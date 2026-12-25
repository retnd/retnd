package state

import (
	"testing"
	"time"
)

func TestIssue1831_TheTimeOfTheLatestBadNewsComesOnlyFromChecksThatWentBad(t *testing.T) {
	failed := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	tested := failed.Add(24 * time.Hour)
	nextDue := failed.Add(90 * 24 * time.Hour)
	for _, c := range []struct {
		name     string
		recovery string
		scrub    *time.Time
		want     time.Time
		bad      bool
	}{
		{"an old scrub failure and a passing recovery test", "passed", &failed, failed, true},
		{"a failed recovery test counts from when it ran", RecoveryFailed, nil, tested, true},
		{"an unfinished recovery test counts from its next try", RecoveryCouldNotComplete, nil, nextDue, true},
		{"nothing bad", "passed", nil, time.Time{}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := Assurance{
				LastFailureAt:     c.scrub,
				RecoveryState:     c.recovery,
				RecoveryTestedAt:  &tested,
				RecoveryNextDueAt: &nextDue,
			}
			at, bad := a.BadNewsAt()
			if bad != c.bad || !at.Equal(c.want) {
				t.Fatalf("got %v %v, want %v %v", at, bad, c.want, c.bad)
			}
		})
	}
}
